package relay

import (
	"bytes"
	"errors"
	"slices"
	"strings"
	"testing"
)

// removalRow is a registrable header removal, as data: E-24's id, one
// removable header of the answer a recipient's gateway relays into the
// network, no inputs, no path, dropping nothing.
func removalRow() Edit {
	return Edit{ID: EditAnswerLocationRemove, Name: "removal", Role: RoleRecipient, Direction: DirectionResponse,
		Kind: EditKindRemoveHeader, Header: "Location"}
}

// A header removal is registrable as one removable header of the answer a
// recipient's gateway relays into the network, with no inputs, at no JSON
// path, dropping no header: its ETag is kept, since the body is not changed.
// Each departure is refused, and only E-24's row may be a removal.
func TestValidateEdits_AHeaderRemoval(t *testing.T) {
	// The headers a removal may remove: a closed list, a reviewed change.
	if got := RemovableHeaders(); !slices.Equal(got, []string{"Location"}) {
		t.Fatalf("RemovableHeaders() = %q, want [Location]", got)
	}
	if err := ValidateEdits([]Edit{removalRow()}); err != nil {
		t.Fatalf("a header removal: %v", err)
	}
	for name, c := range map[string]struct {
		mutate func(*Edit)
		want   string
	}{
		"made on a request":                {func(e *Edit) { e.Direction = DirectionRequest }, "is not made on the answer a recipient's gateway relays"},
		"made by the requester's gateway":  {func(e *Edit) { e.Role = RoleRequester }, "is not made on the answer a recipient's gateway relays"},
		"no header":                        {func(e *Edit) { e.Header = "" }, "not a header a removal may remove"},
		"the listed header misspelled":     {func(e *Edit) { e.Header = "location" }, "not a header a removal may remove"},
		"the ETag":                         {func(e *Edit) { e.Header = "ETag" }, "not a header a removal may remove"},
		"the Content-Type":                 {func(e *Edit) { e.Header = "Content-Type" }, "not a header a removal may remove"},
		"the Retry-After":                  {func(e *Edit) { e.Header = "Retry-After" }, "not a header a removal may remove"},
		"the edit disclosure":              {func(e *Edit) { e.Header = "X-SHN-Edited" }, "not a header a removal may remove"},
		"an input":                         {func(e *Edit) { e.HeaderInputs = []string{TaskLocationInputBase} }, "names inputs"},
		"a JSON path":                      {func(e *Edit) { e.Paths = []string{"$.id"} }, "names a JSON path"},
		"drops the ETag":                   {func(e *Edit) { e.DropsAnswerHeaders = []string{ETagHeader} }, "drops [ETag]"},
		"another id as a removal":          {func(e *Edit) { e.ID = EditCDexTaskLocationRekey }, "a header edit's row, and only one, is of kind set-header"},
		"a body edit's id as a removal":    {func(e *Edit) { e.ID = EditPASPendReturnRekey }, "a header removal's row, and only one, is of kind remove-header"},
		"E-24 as a header edit":            {func(e *Edit) { e.Kind = EditKindSetHeader }, "a header edit's row, and only one, is of kind set-header"},
		"E-24 as a body edit of an answer": {func(e *Edit) { e.Kind = EditKindRemoveMember }, "a header removal's row, and only one, is of kind remove-header"},
	} {
		t.Run(name, func(t *testing.T) {
			row := removalRow()
			c.mutate(&row)
			if err := ValidateEdits([]Edit{row}); err == nil || !strings.Contains(err.Error(), c.want) {
				t.Fatalf("ValidateEdits = %v, want an error containing %q", err, c.want)
			}
		})
	}
}

// HeaderRemoved names the removal on a participant's own answer, relayed
// exactly or body-edited, and keeps every byte of the body and its media
// type; it is refused for anything else: an id that is not a removal or not
// in the registry, a header other than the row's, the gateway's own message,
// transformed or not, a payload that carries a header or query edit, and a
// second removal.
func TestHeaderRemoved(t *testing.T) {
	rows := []Edit{removalRow(), headerRow()}
	body := []byte(`{"resourceType":"Bundle","type":"collection"}`)
	src := Exact(NewBody(body, OriginUpstreamResponse), "application/fhir+json")
	got, err := HeaderRemoved(rows, src, EditAnswerLocationRemove, "location")
	if err != nil {
		t.Fatalf("HeaderRemoved: %v", err)
	}
	if got.Ownership() != OwnershipEdited || !slices.Equal(got.Edits(), []EditID{EditAnswerLocationRemove}) {
		t.Fatalf("ownership %s, edits %v; want edited, [E-24]", got.Ownership(), got.Edits())
	}
	if b := mustTransmit(t, got); !bytes.Equal(b, body) || got.ContentType() != "application/fhir+json" {
		t.Fatalf("the removal changed the body or its media type: %s %q", b, got.ContentType())
	}
	authored, err := Authored(BuilderGatewayRefusal, body, "application/fhir+json")
	if err != nil {
		t.Fatal(err)
	}
	headerEdited, err := HeaderEdited(rows, src, EditCDexTaskLocationRekey, "Location", "https://payer.example/Task/1", toyInputs)
	if err != nil {
		t.Fatal(err)
	}
	queryEdited, err := QueryEdited(Exact(NewBody(nil, OriginPeerFrame), ""), EditSubscriptionURLSearchRekey, "", "url="+addr, e21In)
	if err != nil {
		t.Fatal(err)
	}
	transformed, err := Transformed(authored, EditRegisteredTransform, []byte(`{"a":2}`), func([]byte) ([]byte, error) { return []byte(`{"a":2}`), nil })
	if err != nil {
		t.Fatal(err)
	}
	// A body edit's answer: the removal is made on it too, and names both.
	in := NewBody([]byte(`{"a":1}`), OriginUpstreamResponse)
	d, err := Doc(in)
	if err != nil {
		t.Fatal(err)
	}
	a, _ := d.Member(0, "a")
	bodyEdited, err := Apply(in, "application/json", EditPASPendReturnRekey, d.Replace(a, []byte(`2`)))
	if err != nil {
		t.Fatal(err)
	}
	both, err := HeaderRemoved(rows, bodyEdited, EditAnswerLocationRemove, "Location")
	if err != nil || both.Ownership() != OwnershipEdited || !slices.Equal(both.Edits(), []EditID{EditPASPendReturnRekey, EditAnswerLocationRemove}) {
		t.Fatalf("a body-edited answer: %s %v (%v), want edited by E-10 and E-24", both.Ownership(), both.Edits(), err)
	}
	if b := mustTransmit(t, both); !bytes.Equal(b, mustTransmit(t, bodyEdited)) {
		t.Fatalf("the removal changed the body-edited bytes: %s", b)
	}
	for name, c := range map[string]struct {
		rows   []Edit
		src    Payload
		id     EditID
		header string
		want   error
	}{
		"an id outside the closed set":  {rows, src, "E-99", "Location", ErrUnknownEdit},
		"a removal not in the registry": {[]Edit{headerRow()}, src, EditAnswerLocationRemove, "Location", ErrUnknownEdit},
		"a header edit's id":            {rows, src, EditCDexTaskLocationRekey, "Location", ErrInvalidEdit},
		"another header":                {rows, src, EditAnswerLocationRemove, "ETag", ErrInvalidEdit},
		"the gateway's own message":     {rows, authored, EditAnswerLocationRemove, "Location", ErrInvalidEdit},
		"the zero payload":              {rows, Payload{}, EditAnswerLocationRemove, "Location", ErrInvalidEdit},
		"a header-edited payload":       {rows, headerEdited, EditAnswerLocationRemove, "Location", ErrInvalidEdit},
		"a second removal":              {rows, got, EditAnswerLocationRemove, "Location", ErrInvalidEdit},
		"a query-edited payload":        {rows, queryEdited, EditAnswerLocationRemove, "Location", ErrInvalidEdit},
		"a transformed payload":         {rows, transformed, EditAnswerLocationRemove, "Location", ErrInvalidEdit},
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := HeaderRemoved(c.rows, c.src, c.id, c.header); !errors.Is(err, c.want) {
				t.Fatalf("HeaderRemoved = %v, want %v", err, c.want)
			}
		})
	}
	// A removal is made only by HeaderRemoved, never by ApplyChanges.
	if _, err := ApplyChanges(NewBody(body, OriginUpstreamResponse), "application/fhir+json", Change{Edit: EditAnswerLocationRemove}); !errors.Is(err, ErrInvalidEdit) || !strings.Contains(err.Error(), "made only by HeaderRemoved") {
		t.Fatalf("ApplyChanges with E-24 = %v, want refused", err)
	}
}
