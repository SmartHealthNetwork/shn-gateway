package engine

import (
	"net/http"

	shnsdk "github.com/SmartHealthNetwork/shn-sdk"
)

// backendRequestHeaders are the header fields this gateway sets itself on a
// request to its participant's own system: the credential, the media types,
// the leg's id (CorrelationHeader), the sender the network authenticated
// (RequesterHeader), the edits the network discloses (EditedHeader) and a
// subscriber's own conditions on a call of its Subscription (If-Match,
// Prefer). Each value is the gateway's or the network's statement, so a
// participant's fixed request headers (WithBackendHeaders) may name none of
// them: a configured value would ride on every request where the gateway
// sets none, as if the gateway had stated it. TestBackendRequestHeaders_*
// fails when a request to the participant's system carries a header the
// gateway set that this list does not name.
var backendRequestHeaders = []string{
	"Authorization",
	"Content-Type",
	"Accept",
	CorrelationHeader,
	RequesterHeader,
	EditedHeader,
	shnsdk.FrameHeaderIfMatch,
	shnsdk.FrameHeaderPrefer,
}

// BackendRequestHeaders returns the header fields this gateway sets itself on
// a request to its participant's own system, canonicalized: the names its
// participant's fixed request headers (PAYER_DAVINCI_BACKEND_HEADERS) may not
// set.
func BackendRequestHeaders() []string {
	out := make([]string, len(backendRequestHeaders))
	for i, name := range backendRequestHeaders {
		out[i] = http.CanonicalHeaderKey(name)
	}
	return out
}
