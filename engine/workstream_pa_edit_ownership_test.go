//go:build !shn_coreonly

package engine

import (
	"fmt"
	"maps"
	"slices"
	"strings"
	"testing"

	"github.com/SmartHealthNetwork/shn-gateway/engine/relay"
)

// editTransmit is one transmit an edit is made at: its leg, the role whose
// gateway makes it and the direction of the message it changes.
type editTransmit struct {
	id   relay.EditID
	leg  string
	role relay.Role
	dir  relay.Direction
}

func (t editTransmit) String() string {
	return fmt.Sprintf("%s on %s %s %s", t.id, t.leg, t.role, t.dir)
}

// editOwnershipMismatches compares, edit by edit, the transmits an edit's
// registered row names (its Legs, Role and Direction) with the transmits the
// ownership table permits it at (every key whose rule lists it, as an edit or
// an input edit), and returns each transmit only one of them names, sorted.
// Prime directive 3: every change belongs to a closed, registered set, so an
// edit the table permits where its row does not name it is an edit outside
// that set, and a transmit its row names where the table permits it nowhere
// is a registration the gateway cannot honour.
func editOwnershipMismatches(edits []relay.Edit, table map[relay.Key]relay.Rule) []string {
	registered := map[editTransmit]bool{}
	for _, e := range edits {
		for _, leg := range e.Legs {
			registered[editTransmit{e.ID, leg, e.Role, e.Direction}] = true
		}
	}
	permitted := map[editTransmit]bool{}
	for k, r := range table {
		for _, id := range slices.Concat(r.Edits, r.InputEdits) {
			permitted[editTransmit{id, k.Leg, k.Role, k.Direction}] = true
		}
	}
	var out []string
	for t := range permitted {
		if !registered[t] {
			out = append(out, t.String()+": the ownership table permits it, and its registered row does not name the transmit")
		}
	}
	for t := range registered {
		if !permitted[t] {
			out = append(out, t.String()+": its registered row names the transmit, and no ownership entry permits it")
		}
	}
	slices.Sort(out)
	return out
}

// TestEditOwnershipIsTheRegistry holds, for every registered edit, the
// transmits the ownership table permits it at to be exactly the transmits its
// registered row names: the legs, role and direction of each. It reads the
// gathered registry and the registered table, so it covers every edit of
// every compiled-in workstream.
func TestEditOwnershipIsTheRegistry(t *testing.T) {
	if len(relayEdits) == 0 {
		t.Fatal("fixture: no edits registered")
	}
	for _, m := range editOwnershipMismatches(relayEdits, relay.LegOwnership()) {
		t.Error(m)
	}
	// Every registered edit is permitted somewhere, so no row is left
	// unchecked by having no legs.
	for _, e := range relayEdits {
		if len(e.Legs) == 0 {
			t.Errorf("%s: its registered row names no leg", e.ID)
		}
	}
}

// The guard refuses an ownership entry its edit's registered row does not
// name (on another leg, in another role, in the other direction, and as an
// input edit) and a registered leg no ownership entry permits the edit on.
func TestEditOwnershipGuardRejects(t *testing.T) {
	cloneEdits := func() []relay.Edit {
		out := slices.Clone(relayEdits)
		for i := range out {
			out[i].Legs = slices.Clone(out[i].Legs)
		}
		return out
	}
	withRule := func(k relay.Key, r relay.Rule) map[relay.Key]relay.Rule {
		m := maps.Clone(relay.LegOwnership())
		m[k] = r
		return m
	}
	key := func(leg string, role relay.Role, dir relay.Direction, o relay.Outcome) relay.Key {
		return relay.Key{Leg: leg, Role: role, Direction: dir, Outcome: o}
	}
	removed := relay.Rule{Allowed: []relay.Ownership{relay.OwnershipRelayed, relay.OwnershipEdited}, Edits: []relay.EditID{relay.EditAnswerLocationRemove}}
	e24Leg := cloneEdits()
	for i := range e24Leg {
		if e24Leg[i].ID == relay.EditAnswerLocationRemove {
			e24Leg[i].Legs = append(e24Leg[i].Legs, "cdex-task-status")
		}
	}
	e13Dropped := maps.Clone(relay.LegOwnership())
	k13 := key("cdex-attachment-submit", relay.RoleRecipient, relay.DirectionRequest, relay.OutcomeCarried)
	if r := e13Dropped[k13]; !slices.Contains(r.Edits, relay.EditDTRAdaptiveAddressRestore) {
		t.Fatalf("fixture: %s does not list E-13", k13)
	}
	e13Dropped[k13] = relay.Rule{Allowed: []relay.Ownership{relay.OwnershipRelayed}}
	inputPASClaim := key("pas-claim", relay.RoleRequester, relay.DirectionRequest, relay.OutcomeOriginated)
	inputRule := relay.LegOwnership()[inputPASClaim]
	inputRule.InputEdits = append(slices.Clone(inputRule.InputEdits), relay.EditFacilityReportSubjectRekey)
	for name, c := range map[string]struct {
		edits []relay.Edit
		table map[relay.Key]relay.Rule
		want  string
	}{
		"an ownership entry on a leg its row does not name": {
			relayEdits, withRule(key("cdex-attachment-request", relay.RoleRecipient, relay.DirectionResponse, relay.OutcomeAnswered), removed),
			editTransmit{relay.EditAnswerLocationRemove, "cdex-attachment-request", relay.RoleRecipient, relay.DirectionResponse}.String() + ": the ownership table permits it",
		},
		"an ownership entry on its leg in another role": {
			relayEdits, withRule(key("crd-order-dispatch", relay.RoleRequester, relay.DirectionResponse, relay.OutcomeAnswered), removed),
			editTransmit{relay.EditAnswerLocationRemove, "crd-order-dispatch", relay.RoleRequester, relay.DirectionResponse}.String() + ": the ownership table permits it",
		},
		"an ownership entry on its leg in the other direction": {
			relayEdits, withRule(key("crd-order-dispatch", relay.RoleRecipient, relay.DirectionRequest, relay.OutcomeCarried), removed),
			editTransmit{relay.EditAnswerLocationRemove, "crd-order-dispatch", relay.RoleRecipient, relay.DirectionRequest}.String() + ": the ownership table permits it",
		},
		"an input edit on a leg its row does not name": {
			relayEdits, withRule(inputPASClaim, inputRule),
			editTransmit{relay.EditFacilityReportSubjectRekey, "pas-claim", relay.RoleRequester, relay.DirectionRequest}.String() + ": the ownership table permits it",
		},
		"a registered leg with no ownership entry": {
			e24Leg, relay.LegOwnership(),
			editTransmit{relay.EditAnswerLocationRemove, "cdex-task-status", relay.RoleRecipient, relay.DirectionResponse}.String() + ": its registered row names the transmit, and no ownership entry",
		},
		"a registered leg whose ownership entry no longer lists it": {
			relayEdits, e13Dropped,
			editTransmit{relay.EditDTRAdaptiveAddressRestore, "cdex-attachment-submit", relay.RoleRecipient, relay.DirectionRequest}.String() + ": its registered row names the transmit, and no ownership entry",
		},
	} {
		got := editOwnershipMismatches(c.edits, c.table)
		if !slices.ContainsFunc(got, func(m string) bool { return strings.HasPrefix(m, c.want) }) {
			t.Errorf("%s: mismatches %q, want one starting %q", name, got, c.want)
		}
	}
}
