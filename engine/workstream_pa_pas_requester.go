//go:build !shn_coreonly

package engine

import (
	"context"
	"slices"

	"github.com/SmartHealthNetwork/shn-gateway/internal/pasgraph"
)

// PASRequesterDiffersEvent is the observer event a payer's gateway raises
// when a provider's PAS request (a submission, an update or an inquiry) names
// as its provider an organization none of whose NPIs the network attests for
// the provider that sent it, or names one that cannot be read
// (pasgraph.ClaimProviderNPIs). The request is carried as sent: the payer's
// system, which is told the sender (RequesterHeader) and reads the claim,
// decides what a difference means to it. The event carries no identifier.
// The claim's X12 sender code is not compared: the registry attests none.
const PASRequesterDiffersEvent = "pas.requester-differs"

// notePASRequester raises PASRequesterDiffersEvent for the PAS request bundle
// on leg when its provider organization's NPIs are not the sender's, as the
// leg states the sender (requesterstatement.go). A request that names no
// organization NPI to compare raises nothing.
func (g *Gateway) notePASRequester(ctx context.Context, bundle []byte, corrID, leg string) {
	sender, ok := requesterStatementFrom(ctx)
	if !ok {
		return
	}
	npis, read := pasgraph.ClaimProviderNPIs(bundle)
	differs := read == pasgraph.ProviderUnreadable
	if read == pasgraph.ProviderStated {
		differs = true
		for _, a := range sender.providerIDs {
			if a.System == pasgraph.NPISystem && slices.Contains(npis, a.Value) {
				differs = false
				break
			}
		}
	}
	if differs {
		g.observe(ObserverEvent{Kind: PASRequesterDiffersEvent, Direction: "ingress", LegType: leg, CorrelationID: corrID})
	}
}
