//go:build !shn_coreonly

package engine

import (
	"fmt"
	"strings"

	"github.com/SmartHealthNetwork/shn-gateway/engine/relay"
)

// relayedAnswer is the payer's system's 2xx answer up, relayed into the
// network with media type ct, on a CDS Hooks, DTR, PAS, coverage eligibility
// or CDex attachment submission leg: exactly, or, when the system answered
// with a Location, without it (E-24). The Location names an address in the
// payer's own system, which the provider's system cannot reach through the
// network; the body is the payer's, unchanged, so its ETag is kept. The
// payer's exchange record names the edit (AnswerEdits).
//
// The core refusing the removal is this gateway's fault, never the payer's:
// the error is the leg's no-answer fault (engine 500), so the answer is never
// sent with the Location left out unrecorded. The payload returned with an
// error is HeaderRemoved's zero payload, which no leg admits either.
func relayedAnswer(up upstreamReply, ct string) (relay.Payload, error) {
	p := relay.Exact(up.body, ct)
	if !statesLocation(up.locations) {
		return p, nil
	}
	removed, err := headerRemoved(p, relay.EditAnswerLocationRemove, "Location")
	if err != nil {
		return removed, fmt.Errorf("the answer's Location could not be removed (%s): %w", relay.EditAnswerLocationRemove, err)
	}
	return removed, nil
}

// statesLocation reports whether an answer's Location values state one: a
// value that is not empty once its surrounding whitespace is trimmed.
func statesLocation(values []string) bool {
	for _, v := range values {
		if strings.TrimSpace(v) != "" {
			return true
		}
	}
	return false
}
