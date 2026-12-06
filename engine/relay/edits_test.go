package relay

import (
	"slices"
	"strings"
	"testing"
)

// editRows is one edit per closed id, the rows a registry may hold: a header
// edit's row sets one header of an answer and names the inputs the core's
// check of its id reads.
func editRows() []Edit {
	var rows []Edit
	for _, id := range EditIDs() {
		row := Edit{ID: id, Name: "name-" + string(id), Role: RoleRequester, Direction: DirectionRequest}
		if slices.Contains(headerEdits, id) {
			row.Direction, row.Kind, row.Header, row.HeaderInputs = DirectionResponse, EditKindSetHeader, "Location", headerVerifiers[id].names()
		}
		if slices.Contains(queryEdits, id) {
			row.Role, row.Kind = RoleRecipient, EditKindRewriteQuery
		}
		if slices.Contains(headerRemovals, id) {
			row.Role, row.Direction, row.Kind, row.Header = RoleRecipient, DirectionResponse, EditKindRemoveHeader, "Location"
		}
		rows = append(rows, row)
	}
	return rows
}

// The closed set, once each, is a registry; an id outside the closed set, or
// one two edits declare, is refused.
func TestValidateEditsRows(t *testing.T) {
	if err := ValidateEdits(editRows()); err != nil {
		t.Fatalf("the closed set: %v", err)
	}
	if err := ValidateEdits(nil); err != nil {
		t.Fatalf("no edits: %v", err)
	}
	for name, c := range map[string]struct {
		rows []Edit
		want string
	}{
		"an id outside the closed set": {append(editRows(), Edit{ID: "E-99"}), "E-99 is not in the relay package's closed set"},
		"an id two edits declare":      {append(editRows(), Edit{ID: EditCDSCallbackStrip}), "E-01 is declared twice"},
	} {
		if err := ValidateEdits(c.rows); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: error %v, want one containing %q", name, err, c.want)
		}
	}
}

// The lookups read the rows they are given: a held id has its name and its
// receiving party; an id the rows do not hold has neither.
func TestEditLookupsReadTheRows(t *testing.T) {
	rows := []Edit{
		{ID: EditCDSCallbackStrip, Name: "strip", Role: RoleRequester, Direction: DirectionRequest},
		{ID: EditDTRAdaptiveAddressRestore, Name: "restore", Role: RoleRecipient, Direction: DirectionRequest},
		{ID: EditDTRAnswerLineNames, Name: "names", Role: RoleRecipient, Direction: DirectionResponse},
	}
	for _, c := range []struct {
		id   EditID
		name string
		by   Role
		ok   bool
	}{
		{EditCDSCallbackStrip, "strip", RoleRecipient, true},
		{EditDTRAdaptiveAddressRestore, "restore", 0, true},
		{EditDTRAnswerLineNames, "names", RoleRequester, true},
		{EditCDSPrefetchObtain, "", 0, false},
	} {
		if name, ok := EditName(rows, c.id); name != c.name || ok != c.ok {
			t.Errorf("EditName(%s) = %q %v, want %q %v", c.id, name, ok, c.name, c.ok)
		}
		if by, ok := EditReceivedBy(rows, c.id); by != c.by || ok != c.ok {
			t.Errorf("EditReceivedBy(%s) = %v %v, want %v %v", c.id, by, ok, c.by, c.ok)
		}
	}
	if _, ok := EditName(nil, EditCDSCallbackStrip); ok {
		t.Error("no rows named an edit")
	}
}

// An edit of an answer drops its ETag: the bytes the caller receives are not
// the ones that validator named.
func TestValidateEdits_AnAnswerEditDropsItsETag(t *testing.T) {
	row := Edit{ID: EditPASPendReturnRekey, Direction: DirectionResponse}
	if err := ValidateEdits([]Edit{row}); err == nil || !strings.Contains(err.Error(), "ETag") {
		t.Fatalf("got %v", err)
	}
	row.DropsAnswerHeaders = []string{ETagHeader}
	if err := ValidateEdits([]Edit{row}); err != nil {
		t.Fatal(err)
	}
	if err := ValidateEdits([]Edit{{ID: EditPASPendReturnRekey, Direction: DirectionRequest}}); err != nil {
		t.Fatalf("an edit of a request: %v", err)
	}
	if got := EditDropsAnswerHeaders([]Edit{row}, row.ID); !slices.Equal(got, []string{ETagHeader}) {
		t.Fatalf("EditDropsAnswerHeaders %v", got)
	}
}
