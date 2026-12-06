package relay

import (
	"bytes"
	"errors"
	"fmt"
	"maps"
	"mime"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/SmartHealthNetwork/shn-gateway/engine/relay/internal/splice"
)

var (
	// ErrUnsetOwnership: Transmit was handed a Payload that no constructor
	// made (the zero value, or the result of a refused build).
	ErrUnsetOwnership = errors.New("relay: payload has no ownership")
	// ErrNoOwnershipCheck: Transmit was called without a permission check.
	ErrNoOwnershipCheck = errors.New("relay: transmit needs a permission check")
	// ErrUnknownEdit: Apply names an edit that is not registered, or has no
	// change to apply.
	ErrUnknownEdit = errors.New("relay: unregistered edit")
	// ErrInvalidEdit: an edit operation cannot be applied to the body (a
	// missing or wrong-kind target, an invalid value, overlapping
	// operations, or a name the object already has). This is a fault in the
	// gateway, not in the peer's message.
	ErrInvalidEdit = errors.New("relay: edit cannot be applied")
	// ErrUnknownBuilder: Authored names a builder that is not registered.
	ErrUnknownBuilder = errors.New("relay: unregistered builder")
	// ErrReservedBuilder: Authored names the builder id reserved for tests.
	ErrReservedBuilder = errors.New("relay: reserved builder id")
	// ErrContentType: Authored was given an empty or malformed media type.
	ErrContentType = errors.New("relay: invalid content type")
	// ErrEmbedMismatch: a declared embedded span is not a byte-identical,
	// whole JSON value copied from its source.
	ErrEmbedMismatch = errors.New("relay: embedded span does not match its source")
)

// Ownership says whose message a Payload is. The zero value is invalid.
type Ownership uint8

const (
	// OwnershipRelayed: a peer's message, byte for byte.
	OwnershipRelayed Ownership = iota + 1
	// OwnershipEdited: a peer's message with registered, verified edits.
	OwnershipEdited
	// OwnershipAuthored: the gateway's own message from a registered
	// builder.
	OwnershipAuthored
)

func (o Ownership) String() string {
	switch o {
	case 0:
		return "unset"
	case OwnershipRelayed:
		return "relayed"
	case OwnershipEdited:
		return "edited"
	case OwnershipAuthored:
		return "authored"
	}
	return "Ownership(" + strconv.Itoa(int(o)) + ")"
}

// EditID names a registered edit. The set is closed; each edit is
// disclosed to participants. A retired id is never reused: E-03 (the payer
// identity mapping) is retired, and E-15 was never registered.
type EditID string

const (
	// EditCDSCallbackStrip removes a CDS Hooks request's fhirServer and
	// fhirAuthorization, so a payer never receives a route into the
	// provider's system.
	EditCDSCallbackStrip EditID = "E-01"
	// EditCDSPrefetchObtain adds a prefetch value the request left out,
	// read from the provider's own system.
	EditCDSPrefetchObtain EditID = "E-02"
	// EditDTRCoverageObtain adds the patient's Coverage to a questionnaire
	// package request that carried none, read from the provider's own
	// system.
	EditDTRCoverageObtain EditID = "E-04"
	// EditDTRPatientObtain adds the provider's own Patient record for the bound
	// patient, as a referenced resource, to a questionnaire package request
	// that carried no Patient, so a payer that does not hold the member binds
	// the same subject from the request. An enrichment: not applied to
	// Da Vinci-native traffic unless the participant opts in.
	EditDTRPatientObtain EditID = "E-05"
	// EditEvidenceSubjectRekey re-points the subject.reference of a record a
	// provider's gateway reads from its system of record and puts inside a
	// request it builds (the supplemental report a claim update carries, the
	// evidence a provider-data PAS request carries), from the system's own
	// Patient to the member's network patient, and only when the record names
	// that Patient. An input edit (InputEdited): the request is the builder's
	// own and names it.
	EditEvidenceSubjectRekey EditID = "E-06"
	// EditCDSCoverageCarry carries, as a CDS Hooks request's
	// prefetch.coverage, the Coverage the provider's gateway read through the
	// request's own fhirServer to route by, compensating for the callback
	// strip (EditCDSCallbackStrip), which leaves the payer no way to read it.
	EditCDSCoverageCarry EditID = "E-07"
	// EditDTRAnswerLineNames renames the parameters of a questionnaire
	// package answer whose names belong to another DTR line than the one the
	// requesting participant speaks, to that line's names, so its system finds
	// the package and the outcome under the names its line gives them.
	EditDTRAnswerLineNames EditID = "E-08"
	// EditPASPendReturnRekey re-keys the payer-url input of a PAS Task in a
	// payer's answer, as the provider's gateway relays it to its own
	// system, to the gateway's network return path for the payer that
	// answered, so documentation sent there stays on the network. It is
	// made even where a signature covers the payer-url, and disclosed
	// (signedExempt).
	EditPASPendReturnRekey EditID = "E-10"
	// EditCDexTaskReturnRekey re-keys the payer-url input of a payer's CDex
	// attachment-request Task, as the provider's gateway carries it to its
	// own system, to the gateway's network return path for the payer that
	// sent it, so the documentation the provider sends there stays on the
	// network. It is made even where a signature covers the payer-url, and
	// disclosed (signedExempt).
	EditCDexTaskReturnRekey EditID = "E-11"
	// EditDTRAdaptiveAddressRekey re-keys the questionnaireAdaptive address
	// of each Questionnaire in a questionnaire-fetch answer, as the
	// provider's gateway relays it to its own DTR client, to the gateway's
	// per-payer address for it, so the client's adaptive rounds stay on the
	// network; a boolean true is made explicit as the address. It is made
	// even where a signature covers the address (signedExempt).
	EditDTRAdaptiveAddressRekey EditID = "E-12"
	// EditDTRAdaptiveAddressRestore restores, on a request the payer's
	// gateway forwards to its own system, an address the re-key wrote to the
	// one the payer issued, or to the boolean true, so the payer's system
	// receives the bytes it wrote. It is made even where a signature covers
	// the address (signedExempt).
	EditDTRAdaptiveAddressRestore EditID = "E-13"
	// EditFacilityReportSubjectRekey re-points the subject.reference of a
	// facility's report, read on the federated-query leg, that a provider's
	// gateway puts inside the claim update it builds, to the Claim's patient,
	// once the report is shown to be about that patient; every other byte of
	// the report, the rest of its subject included, is the facility's. An
	// input edit (InputEdited): the update is the builder's own and names it.
	EditFacilityReportSubjectRekey EditID = "E-14"
	// EditCDexTaskLocationRekey writes, on the 2xx answer to a payer's CDex
	// attachment-request Task that the payer's gateway relays to its own
	// system, a Location naming the created Task at the gateway's own base for
	// the provider it was routed to: that base, then the tail the provider's
	// gateway framed from its system's own Location. A header edit
	// (HeaderEdited): no byte of the body changes, so its ETag is kept.
	EditCDexTaskLocationRekey EditID = "E-16"
	// EditSubscriptionEndpointRekey re-keys, on a payer's topic Subscription
	// create or update the provider's gateway forwards to its own system, the
	// Subscription's channel.endpoint to the gateway's own notification
	// address for the subscriber, and its channel.header to exactly two
	// values: the gateway's credential for that address and the subscriber's
	// sealed headers. It is made
	// even where a signature covers the channel, and disclosed, as a signed
	// payer-url's re-key is (signedExempt).
	EditSubscriptionEndpointRekey EditID = "E-19"
	// EditSubscriptionURLSearchRekey re-keys, on a payer's Subscription search
	// the provider's gateway forwards to its own system, the search's url
	// parameter to the notification address EditSubscriptionEndpointRekey
	// would write for the subscriber. A query edit
	// (QueryEdited): no byte of the body changes; the request's query does.
	EditSubscriptionURLSearchRekey EditID = "E-21"
	// EditSubscriptionHeaderSeal seals the channel of a subscriber's topic
	// Subscription create or update its own gateway sends to the network: it
	// removes channel.endpoint and channel.header from the body, and both
	// travel only sealed, in the request frame. It is made even where a signature covers the
	// channel, and
	// disclosed (signedExempt).
	EditSubscriptionHeaderSeal EditID = "E-18"
	// EditSubscriptionEndpointRestore restores, on the notifier's 2xx answer
	// the subscriber's gateway relays to its own system, each Subscription's
	// channel.endpoint and channel.header to what the subscriber wrote, from
	// the sealed values its notification address and X-SHN-Channel header
	// carry, and re-keys each fullUrl and paging link under the notifier's
	// stated base to the subscriber's per-counterpart base. It
	// is made even where a signature covers what it changes, and disclosed
	// (signedExempt).
	EditSubscriptionEndpointRestore EditID = "E-20"
	// EditSubscriptionLocationRekey writes, on the notifier's 2xx answer to a
	// subscriber's Subscription create or update that the subscriber's
	// gateway relays to its own system, a Location naming the Subscription at
	// the gateway's per-counterpart base: that base, then the tail the
	// notifier's gateway framed from its system's own Location
	// (subscriptionLocation). A header edit (HeaderEdited): no byte of the
	// body changes.
	EditSubscriptionLocationRekey EditID = "E-23"
	// EditAnswerLocationRemove removes, from a participant's 2xx answer on a
	// prior-authorization leg that its gateway relays into the network, the
	// Location its system answered with: an address into that system, which
	// the requester cannot reach through the network. A header removal
	// (HeaderRemoved): no byte of the body changes, so its ETag is kept.
	EditAnswerLocationRemove EditID = "E-24"
	// EditCDexTaskNotificationAddressRekey re-keys, on a provider's CDex Task
	// notification the payer's gateway delivers to its own system's
	// notification endpoint, each absolute address into the provider's FHIR
	// server, under the base the provider's gateway stated in the request
	// frame (statedBase), to the payer gateway's own base for that provider:
	// the SubscriptionStatus's subscription and notification-event focus
	// references, each entry.request.url, and each entry.fullUrl that is not a
	// urn:uuid (the payer reads its Task through the
	// network). It is made even where a signature covers what it changes
	// (signedExempt), as E-12 is.
	EditCDexTaskNotificationAddressRekey EditID = "E-17"
	// EditPASNotifiedReturnRekey makes EditPASPendReturnRekey's change on a
	// payer's PAS content notification the provider's gateway delivers to its
	// own system's notification endpoint: each PAS Task's payer-url input in
	// the notified decision re-keyed to the gateway's network return path for
	// the payer that sent it, so documentation sent there stays on the
	// network, as a pended PAS answer's payer-url is re-keyed. It is made even where a
	// signature covers the
	// payer-url, and disclosed (signedExempt).
	EditPASNotifiedReturnRekey EditID = "E-22"
	// EditRegisteredTransform carries a message the gateway built itself (an
	// OwnershipAuthored payload) to the peer's IG line through the registered
	// compatibility steps between the two lines. It rewrites the whole body,
	// is verified by running the steps again (Transformed), and keeps the
	// builder: the result is the builder's message, then this edit.
	EditRegisteredTransform EditID = "E-09"
)

var editIDs = []EditID{EditCDSCallbackStrip, EditCDSPrefetchObtain, EditDTRCoverageObtain, EditDTRPatientObtain, EditEvidenceSubjectRekey, EditCDSCoverageCarry, EditDTRAnswerLineNames, EditRegisteredTransform, EditPASPendReturnRekey, EditCDexTaskReturnRekey, EditDTRAdaptiveAddressRekey, EditDTRAdaptiveAddressRestore, EditFacilityReportSubjectRekey, EditCDexTaskLocationRekey,
	EditCDexTaskNotificationAddressRekey, EditSubscriptionHeaderSeal, EditSubscriptionEndpointRekey, EditSubscriptionEndpointRestore, EditSubscriptionURLSearchRekey, EditPASNotifiedReturnRekey, EditSubscriptionLocationRekey,
	EditAnswerLocationRemove}

// transformEdits are the registered edits made by Transformed, never by
// ApplyChanges: whole-body rewrites of the gateway's own message, each kept
// with its builder.
var transformEdits = []EditID{EditRegisteredTransform}

// headerEdits are the registered edits that set one header of an answer and
// change no byte of its body, made only by HeaderEdited, never by
// ApplyChanges: E-16 and E-23. A registry row of one is an EditKindSetHeader
// row, and only theirs is (ValidateEdits).
var headerEdits = []EditID{EditCDexTaskLocationRekey, EditSubscriptionLocationRekey}

// headerRemovals are the registered edits that remove one header of the
// answer a recipient's gateway relays into the network and change no byte of
// its body, made only by HeaderRemoved, never by ApplyChanges: E-24. A
// registry row of one is an EditKindRemoveHeader row, and only theirs is
// (ValidateEdits).
var headerRemovals = []EditID{EditAnswerLocationRemove}

// queryEdits are the registered edits that rewrite one parameter of the query
// of a request the gateway forwards to its own participant's system, and
// change no byte of the body, made only by QueryEdited, never by ApplyChanges:
// E-21. A registry row of one is an EditKindRewriteQuery row, and only theirs
// is (ValidateEdits).
var queryEdits = []EditID{EditSubscriptionURLSearchRekey}

// inputEdits are the registered edits the gateway makes to a participant's
// record before it puts the record inside a message it builds itself: the
// build is the builder's own message, unmodified after it was built, and
// carries the edited record (InputEdited): E-06, and E-14.
var inputEdits = []EditID{EditEvidenceSubjectRekey, EditFacilityReportSubjectRekey}

// EditIDs returns every registered edit id, in order.
func EditIDs() []EditID { return slices.Clone(editIDs) }

// InputEditIDs returns the registered edits a build may carry a record
// changed by (inputEdits), in order.
func InputEditIDs() []EditID { return slices.Clone(inputEdits) }

// TransformEditIDs returns the registered edits a payload keeps its builder
// through (transformEdits), in order. The SDK publishes the same set as
// shnsdk.BuilderKeepingEdits, for the Audit Plane's bound on a module
// record's builder; the platform's SDK parity suite holds the two equal.
func TransformEditIDs() []EditID { return slices.Clone(transformEdits) }

// Payload is a message a gateway may send. Make one with Exact, Apply,
// ApplyChanges or Authored; read its bytes only through Transmit.
type Payload struct {
	c *sealed
}

// sealed sits behind a pointer so that printing a struct that holds a
// Payload shows an address, never the bytes.
type sealed struct {
	b           sealedBytes
	own         Ownership
	edits       []EditID
	builder     BuilderID
	contentType string
	// inputs are the registered input edits (inputEdits) made to a
	// participant's record the gateway's own build carries (InputEdited).
	inputs []EditID
	// signed names the signatures, by carrier, whose covered content an
	// exempt edit changed (signedExempt).
	signed []string
	// header is the one header a header edit sets (HeaderEdited), nil when
	// the payload sets none.
	header *editedHeader
	// query is the request query a query edit wrote (QueryEdited), nil when
	// the payload rewrites none.
	query *string
}

// editedHeader is the header a header edit sets: its name, as its row writes
// it, and the value the core's check of the edit (headerVerifiers, by its id)
// passed.
type editedHeader struct{ name, value string }

// Ownership reports how the payload was made (0 for the zero Payload).
func (p Payload) Ownership() Ownership {
	if p.c == nil {
		return 0
	}
	return p.c.own
}

// Edits returns a copy of the edits applied, in the order declared; nil
// unless the payload is OwnershipEdited.
func (p Payload) Edits() []EditID {
	if p.c == nil {
		return nil
	}
	return slices.Clone(p.c.edits)
}

// InputEdits returns a copy of the registered input edits made to a
// participant's record that the gateway's own build carries, in the order
// made, each once (InputEdited); nil when the build carries no such record.
// They are not Edits: the build is the builder's message as built.
func (p Payload) InputEdits() []EditID {
	if p.c == nil {
		return nil
	}
	return slices.Clone(p.c.inputs)
}

// SignedEdited names, by carrier (as SignedContentError does), each in-payload
// signature whose covered content an edit exempt from the signed-content
// refusal changed, so the forward can disclose it; nil when none did.
func (p Payload) SignedEdited() []string {
	if p.c == nil {
		return nil
	}
	return slices.Clone(p.c.signed)
}

// EditedHeader returns the header a header edit sets on the answer
// (HeaderEdited): its name, as the edit's row writes it, and its verified
// value. ok is false when the payload sets none. The one answer writer writes
// it, after the answer's own headers.
func (p Payload) EditedHeader() (name, value string, ok bool) {
	if p.c == nil || p.c.header == nil {
		return "", "", false
	}
	return p.c.header.name, p.c.header.value, true
}

// EditedQuery returns the request query a query edit wrote (QueryEdited),
// verified by the core's check of that edit; ok is false when the payload
// rewrites none. The forward that sends the payload sends this query.
func (p Payload) EditedQuery() (query string, ok bool) {
	if p.c == nil || p.c.query == nil {
		return "", false
	}
	return *p.c.query, true
}

// Builder returns the builder id of an OwnershipAuthored payload, and of an
// OwnershipEdited payload Transformed made from one: the builder whose message
// it is, before the edit.
func (p Payload) Builder() BuilderID {
	if p.c == nil {
		return ""
	}
	return p.c.builder
}

// ContentType returns the media type the payload is sent with.
func (p Payload) ContentType() string {
	if p.c == nil {
		return ""
	}
	return p.c.contentType
}

// Len returns the payload's length in bytes.
func (p Payload) Len() int {
	if p.c == nil {
		return 0
	}
	return len(p.c.b.get())
}

// Format prints a summary for every verb; the bytes are never printed.
func (p Payload) Format(f fmt.State, _ rune) {
	if p.c == nil {
		fmt.Fprint(f, "relay.Payload{unset}")
		return
	}
	parts := []string{p.c.own.String()}
	if len(p.c.edits) > 0 {
		ids := make([]string, len(p.c.edits))
		for i, e := range p.c.edits {
			ids[i] = string(e)
		}
		parts = append(parts, "["+strings.Join(ids, ",")+"]")
	}
	if p.c.builder != "" {
		parts = append(parts, string(p.c.builder))
	}
	if p.c.header != nil {
		// The header's name only: its value is an address.
		parts = append(parts, "+"+p.c.header.name)
	}
	if p.c.query != nil {
		// That the query is rewritten only: it names an address.
		parts = append(parts, "+query")
	}
	if p.c.contentType != "" {
		parts = append(parts, p.c.contentType)
	}
	parts = append(parts, strconv.Itoa(len(p.c.b.get()))+" bytes")
	fmt.Fprint(f, "relay.Payload{"+strings.Join(parts, " ")+"}")
}

// Exact relays body unchanged.
func Exact(body Body, contentType string) Payload {
	return Payload{c: &sealed{b: seal(body.bytes()), own: OwnershipRelayed, contentType: contentType}}
}

// Change is one registered edit and the operations that carry it out. The
// operations must come from Doc on the same Body.
type Change struct {
	Edit EditID
	Ops  []Op
	// Restore is E-20's inputs (SubscriptionRestoreInputs): the search the
	// subscriber's gateway framed, which the core's check of a restored
	// link's url reads. Only an E-20 change carries it, and only one change
	// of a set; nil is an E-20 change on an answer to no framed search.
	Restore *SubscriptionRestoreInputs
}

// Apply applies one registered edit to body. See ApplyChanges.
func Apply(body Body, contentType string, id EditID, ops ...Op) (Payload, error) {
	return ApplyChanges(body, contentType, Change{Edit: id, Ops: ops})
}

// spliceHook performs the splice; tests replace it to inject faults.
var spliceHook = func(d *splice.Doc, ops ...splice.Op) ([]byte, []splice.Edit, error) {
	return d.Apply(ops...)
}

// ApplyChanges applies registered edits to body, all resolved against the
// body as received, and returns the result as OwnershipEdited.
//
// The body is scanned strictly first (the scan refusals Decode lists). The
// edited bytes are then checked independently of the code that produced them (see
// model.check), and any disagreement is ErrVerifyMismatch:
//
//   - the output is the original with only the splice's reported spans
//     substituted;
//   - each reported span is either exactly a replaced value, or holds at
//     least one declared removal or addition and otherwise only whitespace
//     and commas;
//   - a fresh scan of the output holds exactly the declared values at the
//     declared places, every surviving member keeps its name token byte for
//     byte, and every value no operation addresses is unchanged.
//
// Not pinned byte for byte: the whitespace and the one comma that separate
// a removed or added member (or element) from its neighbours, the spelling
// of an inserted member's name (it is compared after unescaping), and the
// whitespace inside an object the change creates.
//
// A change that would alter content covered by an in-payload signature is
// refused with a *SignedContentError naming the change's edit, except the
// one place an exempt edit may change there (signedExempt): that change is
// made, and SignedEdited names the signatures it covered. An
// operation that leaves the bytes as they were (a same-value replace, or
// ensuring an object that already exists) is not an edit: when no
// operation changes anything, the result is the body relayed exactly, and
// Edits lists only the changes that altered bytes.
func ApplyChanges(body Body, contentType string, changes ...Change) (Payload, error) {
	if len(changes) == 0 {
		return Payload{}, fmt.Errorf("%w: no change given", ErrUnknownEdit)
	}
	for _, c := range changes {
		if !slices.Contains(editIDs, c.Edit) {
			return Payload{}, fmt.Errorf("%w: %q", ErrUnknownEdit, c.Edit)
		}
		if slices.Contains(transformEdits, c.Edit) {
			return Payload{}, fmt.Errorf("%w: %s is made only by Transformed", ErrInvalidEdit, c.Edit)
		}
		if slices.Contains(headerEdits, c.Edit) {
			return Payload{}, fmt.Errorf("%w: %s is made only by HeaderEdited", ErrInvalidEdit, c.Edit)
		}
		if slices.Contains(headerRemovals, c.Edit) {
			return Payload{}, fmt.Errorf("%w: %s is made only by HeaderRemoved", ErrInvalidEdit, c.Edit)
		}
		if slices.Contains(queryEdits, c.Edit) {
			return Payload{}, fmt.Errorf("%w: %s is made only by QueryEdited", ErrInvalidEdit, c.Edit)
		}
	}
	var restoreIn *SubscriptionRestoreInputs
	for _, c := range changes {
		switch {
		case c.Restore == nil:
		case c.Edit != EditSubscriptionEndpointRestore:
			return Payload{}, fmt.Errorf("%w: %s takes no restore inputs; only %s does", ErrInvalidEdit, c.Edit, EditSubscriptionEndpointRestore)
		case restoreIn != nil:
			return Payload{}, fmt.Errorf("%w: two changes carry restore inputs", ErrInvalidEdit)
		default:
			in := *c.Restore
			in.Sealed = slices.Clone(c.Restore.Sealed)
			restoreIn = &in
		}
	}
	src := body.bytes()
	doc, err := scan(src)
	if err != nil {
		return Payload{}, err
	}
	var ops []splice.Op
	for _, c := range changes {
		for _, op := range c.Ops {
			if op.op == nil {
				return Payload{}, fmt.Errorf("%w: zero operation in %s", ErrInvalidEdit, c.Edit)
			}
			if op.body != body.c {
				return Payload{}, fmt.Errorf("%w: an operation in %s was made from another body's Document", ErrInvalidEdit, c.Edit)
			}
			ops = append(ops, op.op)
		}
	}
	// The expected result is derived from the operations before the splice
	// runs, so a faulty splice cannot influence it.
	m, err := buildModel(doc, src, ops)
	if err != nil {
		return Payload{}, fmt.Errorf("%w: %v", ErrInvalidEdit, err)
	}
	m.restoreIn = restoreIn
	out, spans, err := spliceHook(doc, ops...)
	if err != nil {
		// The splice's own errors are reported as text only: a name
		// collision here is the gateway's fault, not a duplicate in the
		// peer's message.
		return Payload{}, fmt.Errorf("%w: %v", ErrInvalidEdit, err)
	}
	if err := m.check(out, spans); err != nil {
		return Payload{}, err
	}
	if bytes.Equal(out, src) {
		return Exact(body, contentType), nil
	}
	cov := coverage(src)
	var applied []EditID
	var signed []string
	inSigned := map[string]bool{} // signed's carriers, so many carriers cost no more than their number
	i := 0
	for _, c := range changes {
		changed := false
		for range c.Ops {
			eff := m.effects[i]
			i++
			if eff == nil {
				continue
			}
			changed = true
			if adaptiveEdits[c.Edit] {
				if err := m.adaptiveChange(c.Edit, *eff); err != nil {
					return Payload{}, err
				}
			}
			carriers := cov.hits(*eff)
			if len(carriers) == 0 {
				continue
			}
			if !m.signedExemption(c.Edit, *eff) {
				return Payload{}, &SignedContentError{Edit: c.Edit, Carrier: carriers[0]}
			}
			for _, carrier := range carriers {
				if !inSigned[carrier] {
					inSigned[carrier] = true
					signed = append(signed, carrier)
				}
			}
		}
		if changed && !slices.Contains(applied, c.Edit) {
			applied = append(applied, c.Edit)
		}
	}
	// After each adaptive edit's own change is checked: over the whole
	// document, no address is added, removed or changed in form but by those.
	if err := m.adaptiveFormsHeld(out, changes); err != nil {
		return Payload{}, err
	}
	// Then an edit with a registered check of its own (bodyEditChecks) is
	// held to it on every change, signed content or not.
	i = 0
	for _, c := range changes {
		for range c.Ops {
			eff := m.effects[i]
			i++
			if check, ok := bodyEditChecks[c.Edit]; ok && eff != nil && !check(m, *eff) {
				return Payload{}, fmt.Errorf("%w: %s changes a place, or writes a value, its registered check does not allow", ErrVerifyMismatch, c.Edit)
			}
		}
	}
	if len(applied) == 0 {
		// The output changed although no operation declares a change.
		return Payload{}, fmt.Errorf("%w: output changed but no operation did", ErrVerifyMismatch)
	}
	return Payload{c: &sealed{b: seal(out), own: OwnershipEdited, edits: applied, contentType: contentType, signed: signed}}, nil
}

// Transformed seals out as src, a message the gateway built (OwnershipAuthored),
// carried through the registered transform id: OwnershipEdited, with id as its
// one edit and src's builder kept.
//
// rederive is the registered steps the transform names, run over src's bytes.
// out is checked against them, independently of the code that produced it:
// rederive runs twice, and both runs must equal out byte for byte. A
// difference between the runs is a step that is not deterministic, and a
// difference from out is output the steps did not make; either is
// ErrVerifyMismatch. src that is not OwnershipAuthored, or an id that is not a
// registered transform, is ErrInvalidEdit (ErrUnknownEdit for an id that is
// not registered at all). When out equals src's bytes no edit was made: src is
// returned and the steps are not run. Otherwise a JSON body out must be one
// well-formed document (see Decode).
func Transformed(src Payload, id EditID, out []byte, rederive func([]byte) ([]byte, error)) (Payload, error) {
	switch {
	case !slices.Contains(editIDs, id):
		return Payload{}, fmt.Errorf("%w: %q", ErrUnknownEdit, id)
	case !slices.Contains(transformEdits, id):
		return Payload{}, fmt.Errorf("%w: %s is not a registered transform", ErrInvalidEdit, id)
	case src.Ownership() != OwnershipAuthored:
		return Payload{}, fmt.Errorf("%w: %s transforms only the gateway's own message, not %s", ErrInvalidEdit, id, src.Ownership())
	case rederive == nil:
		return Payload{}, fmt.Errorf("%w: %s names no steps to verify it against", ErrInvalidEdit, id)
	}
	in := src.c.b.get()
	if bytes.Equal(out, in) {
		return src, nil
	}
	first, err := rederive(bytes.Clone(in))
	if err != nil {
		return Payload{}, fmt.Errorf("%w: %s: the registered steps refused: %v", ErrVerifyMismatch, id, err)
	}
	second, err := rederive(bytes.Clone(in))
	if err != nil {
		return Payload{}, fmt.Errorf("%w: %s: the registered steps refused on a second run: %v", ErrVerifyMismatch, id, err)
	}
	if !bytes.Equal(first, second) {
		return Payload{}, fmt.Errorf("%w: %s: the registered steps are not deterministic", ErrVerifyMismatch, id)
	}
	if !bytes.Equal(first, out) {
		return Payload{}, fmt.Errorf("%w: %s: the output is not what the registered steps make", ErrVerifyMismatch, id)
	}
	if mt, _, err := mime.ParseMediaType(src.c.contentType); err == nil && (mt == "application/json" || strings.HasSuffix(mt, "+json")) && len(out) > 0 {
		if _, err := scan(out); err != nil {
			return Payload{}, err
		}
	}
	return Payload{c: &sealed{b: seal(bytes.Clone(out)), own: OwnershipEdited, edits: []EditID{id}, builder: src.c.builder, contentType: src.c.contentType, inputs: slices.Clone(src.c.inputs)}}, nil
}

// HeaderEdited returns src, a peer's message relayed exactly
// (OwnershipRelayed) or with registered body edits made to it
// (OwnershipEdited by ApplyChanges or Then), with the registered header edit
// id made: OwnershipEdited, with src's edits, then id, src's sealed bytes,
// media type and the signatures its body edits changed (SignedEdited)
// unchanged, and the header id's row names set to value (EditedHeader). A
// header edit changes no byte of the body, so it changes no signed content:
// the signatures src names are its body edits', never id's.
//
// rows is the gateway's registry of edits (ValidateEdits), from which id's row
// is read and checked again (a header edit the core checks, setting a listed
// header). in are the facts value was made from, by the names the row
// declares, all of them and no other. The core decides what the edit touches,
// one listed header and no byte of the body, and checks value with its own
// check of id (headerVerifiers) against in: no row and no caller supplies one.
// value must first be a non-empty HTTP field value a frame and a response can
// carry exactly. Refused: an id that is not registered, in the closed set or
// in rows (ErrUnknownEdit); a row that is not a valid header edit, a header
// other than the row's (compared case-insensitively, as HTTP field names are),
// inputs other than the row's, src that is not relayed exactly, or a value
// that is empty or cannot be carried (ErrInvalidEdit); and a value the core's
// check refuses (ErrVerifyMismatch). An edited src is refused (ErrInvalidEdit)
// when it already carries a header edit, a query edit or a builder (the
// gateway's own message, transformed): a header edit is made once, last, on a
// peer's body.
func HeaderEdited(rows []Edit, src Payload, id EditID, header, value string, in HeaderInputs) (Payload, error) {
	if !slices.Contains(editIDs, id) {
		return Payload{}, fmt.Errorf("%w: %q", ErrUnknownEdit, id)
	}
	row, ok := editIn(rows, id)
	if !ok {
		return Payload{}, fmt.Errorf("%w: %s is not in the registry", ErrUnknownEdit, id)
	}
	if err := validateHeaderEdit(row); err != nil {
		return Payload{}, fmt.Errorf("%w: %v", ErrInvalidEdit, err)
	}
	switch {
	case !strings.EqualFold(header, row.Header):
		return Payload{}, fmt.Errorf("%w: %s sets %s, not %q", ErrInvalidEdit, id, row.Header, header)
	case !sameInputs(in, row.HeaderInputs):
		return Payload{}, fmt.Errorf("%w: %s is made from %v, not the inputs given", ErrInvalidEdit, id, row.HeaderInputs)
	case src.Ownership() != OwnershipRelayed && src.Ownership() != OwnershipEdited:
		return Payload{}, fmt.Errorf("%w: %s is made only on a peer's message, relayed exactly or body-edited, not %s", ErrInvalidEdit, id, src.Ownership())
	case src.c.header != nil || src.c.query != nil || src.c.builder != "":
		return Payload{}, fmt.Errorf("%w: %s is made only on a peer's body, relayed exactly or with body edits alone", ErrInvalidEdit, id)
	case !fieldValue(value):
		return Payload{}, fmt.Errorf("%w: %s: the value is empty or not an HTTP field value", ErrInvalidEdit, id)
	}
	if err := headerVerifiers[id].verify(value, maps.Clone(in)); err != nil {
		return Payload{}, fmt.Errorf("%w: %s: the registered verifier refused the value: %v", ErrVerifyMismatch, id, err)
	}
	edits := append(slices.Clone(src.c.edits), id)
	return Payload{c: &sealed{b: src.c.b, own: OwnershipEdited, edits: edits, contentType: src.c.contentType,
		signed: slices.Clone(src.c.signed), header: &editedHeader{name: row.Header, value: value}}}, nil
}

// HeaderRemoved returns src, its body unchanged, with the header id's row
// names removed from the answer its system gave (a header removal,
// EditKindRemoveHeader): the bytes are src's, and the edit is named on the
// payload, so the answer's record names it. A removal changes no byte of the
// body, so it changes no signed content and keeps the answer's ETag.
//
// rows is the gateway's registry of edits (ValidateEdits), from which id's
// row is read and checked again. Refused: an id that is not registered, in
// the closed set or in rows (ErrUnknownEdit); a row that is not a valid
// header removal, a header other than the row's (compared
// case-insensitively, as HTTP field names are), and src that is not a peer's
// message relayed exactly or body-edited, that carries a header edit, a
// query edit or a builder, or that already names id (ErrInvalidEdit): a
// removal is made once, on a participant's own answer.
func HeaderRemoved(rows []Edit, src Payload, id EditID, header string) (Payload, error) {
	if !slices.Contains(editIDs, id) {
		return Payload{}, fmt.Errorf("%w: %q", ErrUnknownEdit, id)
	}
	row, ok := editIn(rows, id)
	if !ok {
		return Payload{}, fmt.Errorf("%w: %s is not in the registry", ErrUnknownEdit, id)
	}
	if err := validateHeaderRemoval(row); err != nil {
		return Payload{}, fmt.Errorf("%w: %v", ErrInvalidEdit, err)
	}
	switch {
	case !strings.EqualFold(header, row.Header):
		return Payload{}, fmt.Errorf("%w: %s removes %s, not %q", ErrInvalidEdit, id, row.Header, header)
	case src.Ownership() != OwnershipRelayed && src.Ownership() != OwnershipEdited:
		return Payload{}, fmt.Errorf("%w: %s is made only on a peer's message, relayed exactly or body-edited, not %s", ErrInvalidEdit, id, src.Ownership())
	case src.c.header != nil || src.c.query != nil || src.c.builder != "":
		return Payload{}, fmt.Errorf("%w: %s is made only on a peer's body, relayed exactly or with body edits alone", ErrInvalidEdit, id)
	case slices.Contains(src.c.edits, id):
		return Payload{}, fmt.Errorf("%w: %s is made once", ErrInvalidEdit, id)
	}
	edits := append(slices.Clone(src.c.edits), id)
	return Payload{c: &sealed{b: src.c.b, own: OwnershipEdited, edits: edits, contentType: src.c.contentType,
		signed: slices.Clone(src.c.signed), inputs: slices.Clone(src.c.inputs)}}, nil
}

// sameInputs reports whether in names exactly the inputs names declares.
func sameInputs(in HeaderInputs, names []string) bool {
	if len(in) != len(names) {
		return false
	}
	for _, n := range names {
		if _, ok := in[n]; !ok {
			return false
		}
	}
	return true
}

// fieldValue reports whether s is a non-empty HTTP field value a response and
// a frame carry exactly: valid UTF-8, no control character (a horizontal tab
// within it aside) and no space or tab at either end (RFC 9110 section 5.5).
func fieldValue(s string) bool {
	if s == "" || !utf8.ValidString(s) {
		return false
	}
	if c := s[0]; c == ' ' || c == '\t' {
		return false
	}
	if c := s[len(s)-1]; c == ' ' || c == '\t' {
		return false
	}
	for i := 0; i < len(s); i++ {
		if c := s[i]; (c < 0x20 && c != '\t') || c == 0x7f {
			return false
		}
	}
	return true
}

// InputEdited returns src, a message the gateway built (OwnershipAuthored),
// noting that the build carries a participant's record the registered input
// edits ids changed before it was built (E-06: an evidence record read from
// the participant's own system, its subject re-pointed to the member; E-14: a
// facility's report, its subject.reference re-pointed to the Claim's
// patient). The
// result is still OwnershipAuthored under src's builder, with src's bytes:
// the message is the builder's own, unmodified after the build. It names the
// ids in InputEdits, after any src already names, each once, and Transformed
// keeps them.
//
// An id that is not registered is ErrUnknownEdit; one that is not an input
// edit, or src that is not OwnershipAuthored, is ErrInvalidEdit. With no ids,
// src is returned.
func InputEdited(src Payload, ids ...EditID) (Payload, error) {
	for _, id := range ids {
		switch {
		case !slices.Contains(editIDs, id):
			return Payload{}, fmt.Errorf("%w: %q", ErrUnknownEdit, id)
		case !slices.Contains(inputEdits, id):
			return Payload{}, fmt.Errorf("%w: %s is not made to a record a build carries", ErrInvalidEdit, id)
		}
	}
	if src.Ownership() != OwnershipAuthored {
		return Payload{}, fmt.Errorf("%w: input edits are noted only on the gateway's own message, not %s", ErrInvalidEdit, src.Ownership())
	}
	if len(ids) == 0 {
		return src, nil
	}
	c := *src.c
	c.inputs = slices.Clone(src.c.inputs)
	for _, id := range ids {
		if !slices.Contains(c.inputs, id) {
			c.inputs = append(c.inputs, id)
		}
	}
	return Payload{c: &c}, nil
}

// Embed declares that b[At:At+(End-Start)] is a copy of Source's bytes
// [Start, End), which must be one whole JSON value in Source.
type Embed struct {
	Source     Body
	Start, End int
	At         int
}

// Authored seals b as the gateway's own message from builder id.
//
// id must be registered (ErrUnknownBuilder); the id reserved for tests is
// refused (ErrReservedBuilder). contentType must be a valid media type
// (ErrContentType). A non-empty body with a JSON media type
// (application/json or any +json type) must be one well-formed document
// with no repeated member names (see Decode); other media types and empty
// bodies are not scanned. Each embed is verified exactly
// (ErrEmbedMismatch): the source span is a whole JSON value in its source,
// the bytes at At are identical to it, and, when b was scanned, the
// destination is a whole JSON value in b.
func Authored(id BuilderID, b []byte, contentType string, embeds ...Embed) (Payload, error) {
	if id == builderTestInjected {
		return Payload{}, fmt.Errorf("%w: %q", ErrReservedBuilder, id)
	}
	if _, ok := authoredBuilders[id]; !ok {
		return Payload{}, fmt.Errorf("%w: %q", ErrUnknownBuilder, id)
	}
	mt, _, err := mime.ParseMediaType(contentType)
	if err != nil {
		return Payload{}, fmt.Errorf("%w: %q: %v", ErrContentType, contentType, err)
	}
	b = bytes.Clone(b)
	var doc *splice.Doc
	if len(b) > 0 && (mt == "application/json" || strings.HasSuffix(mt, "+json")) {
		if doc, err = scan(b); err != nil {
			return Payload{}, err
		}
	}
	if err := verifyEmbeds(b, doc, embeds); err != nil {
		return Payload{}, err
	}
	return Payload{c: &sealed{b: seal(b), own: OwnershipAuthored, builder: id, contentType: contentType}}, nil
}

// valueSpans maps the start offset of every value in d to its end.
func valueSpans(d *splice.Doc) map[int]int {
	m := make(map[int]int, d.Len())
	for i := 0; i < d.Len(); i++ {
		s, e := d.Span(splice.NodeID(i))
		m[s] = e
	}
	return m
}

// verifyEmbeds checks every embed, scanning each distinct source once.
func verifyEmbeds(b []byte, doc *splice.Doc, embeds []Embed) error {
	if len(embeds) == 0 {
		return nil
	}
	var dst map[int]int
	if doc != nil {
		dst = valueSpans(doc)
	}
	type source struct {
		spans map[int]int
		err   error
	}
	sources := map[*bodyContent]*source{}
	for i, e := range embeds {
		src := sources[e.Source.c]
		if src == nil {
			src = &source{}
			if d, err := scan(e.Source.bytes()); err != nil {
				src.err = err
			} else {
				src.spans = valueSpans(d)
			}
			sources[e.Source.c] = src
		}
		if err := verifyEmbed(b, dst, e, src.spans, src.err); err != nil {
			return fmt.Errorf("%w: embed %d: %v", ErrEmbedMismatch, i, err)
		}
	}
	return nil
}

func verifyEmbed(b []byte, dst map[int]int, e Embed, srcSpans map[int]int, srcErr error) error {
	src := e.Source.bytes()
	if e.Start < 0 || e.End > len(src) || e.Start >= e.End {
		return fmt.Errorf("source span [%d,%d) outside a %d-byte source", e.Start, e.End, len(src))
	}
	n := e.End - e.Start
	if e.At < 0 || e.At > len(b)-n {
		return fmt.Errorf("destination %d+%d outside a %d-byte body", e.At, n, len(b))
	}
	if !bytes.Equal(b[e.At:e.At+n], src[e.Start:e.End]) {
		return fmt.Errorf("bytes at %d differ from the source span", e.At)
	}
	if srcErr != nil {
		return fmt.Errorf("source: %v", srcErr)
	}
	if end, ok := srcSpans[e.Start]; !ok || end != e.End {
		return fmt.Errorf("source span [%d,%d) is not a whole JSON value", e.Start, e.End)
	}
	if dst != nil {
		if end, ok := dst[e.At]; !ok || end != e.At+n {
			return fmt.Errorf("destination [%d,%d) is not a whole JSON value", e.At, e.At+n)
		}
	}
	return nil
}

// Transmit returns a copy of p's bytes for sending, after check admits p.
// A Payload that no constructor made is refused with ErrUnsetOwnership
// before check runs; a nil check is ErrNoOwnershipCheck; a refusal from
// check is returned wrapped. This is the only way to read a Payload's
// bytes.
func Transmit(p Payload, check func(Payload) error) ([]byte, error) {
	if p.Ownership() == 0 {
		return nil, ErrUnsetOwnership
	}
	if check == nil {
		return nil, ErrNoOwnershipCheck
	}
	if err := check(p); err != nil {
		return nil, fmt.Errorf("relay: transmit refused (%s): %w", p.Ownership(), err)
	}
	return bytes.Clone(p.c.b.get()), nil
}
