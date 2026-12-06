package engine

import (
	"context"
	"net/http"
	"slices"
	"strings"

	"github.com/SmartHealthNetwork/shn-gateway/internal/fhirclient"
	shnsdk "github.com/SmartHealthNetwork/shn-sdk"
)

// The requester statement: on a leg that states its requester
// (legSpec.StatesRequester), the recipient's gateway names the participant
// the network authenticated as the leg's sender to its own participant's
// system, on every call it makes there within the leg, in RequesterHeader:
// the sender's participant id, then the identifiers the network's registry
// attests for it. It is the gateway's own statement, from the envelope's
// authenticated sender and the registry, never read from a caller and never
// a change to the sender's message; the participant's system need not read
// it, and nothing the network decides rests on its reading it.
//
// The statement is made only when the network can make it. The inbound route
// refuses a sender its registry does not hold before any leg opens
// (requesterKnown), so the sender's entry is held when the leg opens:
//   - an entry of a role the leg's row takes as its sender's is stated, its
//     attested identifiers listed, or left out when it attests none;
//   - an entry gone by then (dropped mid-leg) states nothing: the leg fails
//     as this gateway's own fault, 500, and nothing is sent, as an answer to
//     such a requester could not be sealed in any case;
//   - an entry of another role does not take the leg: refused 403 on
//     per-leg authority, at every conformance level, with nothing sent. It is
//     reached only where this gateway's registry and the Authorization
//     Framework that minted the leg's token disagree about the sender.
//
// So "attests none" is never stated for a sender the gateway could not read.

// RequesterHeader names, on every call a gateway makes to its participant's
// own system within a leg that states its requester (legSpec.StatesRequester),
// the participant the network authenticated as the leg's sender: its
// participant id, then `; identifiers="<system>|<value> …"`, the identifiers
// the network's registry attests for it, space-separated, when it has any.
// On a payer's attachment request it names the payer that sent the Task, so a
// provider's release decision need not rest on the Task's own requester; on a
// provider's request to a payer (a CRD hook, PAS, eligibility, DTR's
// questionnaire requests, a documentation submission), the provider that sent
// it. The read of a payer's CDS service listing serves every CRD leg rather
// than the one that started it, and names no one. The gateway sets it alone
// and never reads it from a caller.
const RequesterHeader = "X-SHN-Requester"

// requesterStatement is the leg's authenticated sender as its recipient's
// gateway states it: its participant id and the identifiers the registry
// attests for it in its role, a provider's organization identifiers or a
// payer's identities, kept as their own types.
type requesterStatement struct {
	id          string
	providerIDs []shnsdk.ProviderIdentifier
	payerIDs    []shnsdk.PayerIdentifier
}

// header is RequesterHeader's value for s.
func (s requesterStatement) header() string {
	pairs := make([]identifierPair, 0, len(s.providerIDs)+len(s.payerIDs))
	for _, id := range s.providerIDs {
		pairs = append(pairs, identifierPair{id.System, id.Value})
	}
	for _, id := range s.payerIDs {
		pairs = append(pairs, identifierPair{id.System, id.Value})
	}
	return requesterHeaderValue(s.id, pairs)
}

// identifierPair is one attested identifier as RequesterHeader lists it:
// its system and value. The registry's provider and payer identifiers stay
// distinct types (shnsdk.ProviderIdentifier, shnsdk.PayerIdentifier), so one
// is never read as the other; they meet only here, as the header's grammar.
type identifierPair struct{ system, value string }

// requesterHeaderValue is RequesterHeader's value for participant and the
// identifiers the network attests for it: the participant's id, then
// `; identifiers="<system>|<value> …"`, space-separated, when it has any. A
// registry identifier holds no whitespace and no '|' (the registrar's rule),
// so the list reads back unambiguously; a quote or a backslash in one is
// escaped as a quoted-string's.
func requesterHeaderValue(participant string, ids []identifierPair) string {
	if len(ids) == 0 {
		return participant
	}
	parts := make([]string, len(ids))
	for i, id := range ids {
		parts[i] = id.system + "|" + id.value
	}
	esc := strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(strings.Join(parts, " "))
	return participant + `; identifiers="` + esc + `"`
}

// The answers to a sender the network cannot state.
const (
	// errRequesterDropped: the sender's entry left this gateway's registry
	// after the inbound route resolved it.
	errRequesterDropped = "the gateway cannot name the request's sender to its participant's system: the sender left its registry after the request reached it; nothing was sent"
	// errRequesterRole: the sender's registered role is not one the leg takes
	// as its sender's.
	errRequesterRole = "the request's sender is not registered in a role that sends this request; nothing was sent"
)

// stateRequester is the statement of sender on a leg whose row takes roles
// as its sender's. A sender it cannot state is answered: status is 500 for an
// entry not held, this gateway's own fault, or 403 for an entry of
// another role, refused on per-leg authority; msg says which.
func (g *Gateway) stateRequester(sender string, roles []string) (s requesterStatement, status int, msg string) {
	e, ok := g.cfg.Reg.Lookup(sender)
	if !ok {
		return requesterStatement{}, http.StatusInternalServerError, errRequesterDropped
	}
	if !slices.Contains(roles, e.Role) {
		return requesterStatement{}, http.StatusForbidden, errRequesterRole
	}
	s.id = sender
	switch e.Role {
	case "provider":
		s.providerIDs = append([]shnsdk.ProviderIdentifier(nil), e.ProviderIDs...)
	case "payer":
		s.payerIDs = append([]shnsdk.PayerIdentifier(nil), e.PayerIDs...)
	}
	return s, 0, ""
}

type requesterStatementKey struct{}

// withRequesterStatement returns ctx carrying s for every call to this
// gateway's participant's system within the leg: each forward
// (nativeResponder.sendVia) and, on a payer's gateway, each read of its
// system of record (fhirclient.Do), whose answers decide a provider's request
// as the forward's do.
func (g *Gateway) withRequesterStatement(ctx context.Context, s requesterStatement) context.Context {
	ctx = context.WithValue(ctx, requesterStatementKey{}, s)
	if g.cfg.Role == "payer" {
		ctx = fhirclient.WithRequester(ctx, s.header())
	}
	return ctx
}

// requesterStatementFrom is the statement the leg carries; ok is false on a
// leg that states none.
func requesterStatementFrom(ctx context.Context) (requesterStatement, bool) {
	s, ok := ctx.Value(requesterStatementKey{}).(requesterStatement)
	return s, ok
}
