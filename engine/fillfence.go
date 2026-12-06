package engine

import (
	"context"
	"errors"
	"net/http"

	vocab "github.com/SmartHealthNetwork/shn-gateway/recording"
)

// The fill fence's refusals: this gateway never inserts, into a request it
// carries, a record it read that is not the bound patient's own. That is SHN's
// own edit to the message, so it refuses at every level.
const (
	fillFencedBinary       = "system of record returned a Binary resource"
	fillFencedOtherPatient = "system of record returned another patient's resource"
)

// isFillFenced reports whether msg is a fill fence's refusal.
func isFillFenced(msg string) bool {
	return msg == fillFencedBinary || msg == fillFencedOtherPatient
}

// recordAnotherPatients records the refusal of a record the participant's own
// system answered for another patient (a fill fence's, or the fhirServer
// read's) by what it is. A record the gateway adds to the request (added: an
// enrichment's fill, or the fhirServer read's Coverage E-07 carries) is the
// fidelity of this gateway's own edit, refused at its build: a filled value
// is only ever the patient's own, read from the participant's system. One
// read only to route the request by is added to nothing, so no network rule
// refuses it: the participant's own system answered wrongly, and this gateway
// answers for that failure (ExchangeUpstreamError).
func recordAnotherPatients(ctx context.Context, added bool) {
	if added {
		exchangeOf(ctx).refusingFidelity(vocab.RefusalStageBuild)
		return
	}
	exchangeOf(ctx).decided(ExchangeUpstreamError, "", "")
}

// fillFenceRefusal is the refusal for a record the fill fence refused.
func fillFenceRefusal(err error) (int, string) {
	var ce *CompartmentError
	if errors.As(err, &ce) && ce.Reason == opaqueContentReason {
		return http.StatusBadGateway, fillFencedBinary
	}
	return http.StatusBadGateway, fillFencedOtherPatient
}
