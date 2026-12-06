package engine

import (
	"net/http"
	"slices"
	"testing"

	shnsdk "github.com/SmartHealthNetwork/shn-sdk"
)

// The list holds the headers named for what the gateway states: the sender,
// the disclosed edits, the leg's id and the credential, each canonical.
func TestBackendRequestHeaders_NamesTheGatewaysOwnStatements(t *testing.T) {
	listed := BackendRequestHeaders()
	for _, name := range []string{RequesterHeader, EditedHeader, CorrelationHeader, "Authorization", shnsdk.FrameHeaderIfMatch, shnsdk.FrameHeaderPrefer} {
		if !slices.Contains(listed, http.CanonicalHeaderKey(name)) {
			t.Errorf("BackendRequestHeaders does not list %s", name)
		}
	}
	for _, name := range listed {
		if name != http.CanonicalHeaderKey(name) {
			t.Errorf("BackendRequestHeaders lists %q, not canonical", name)
		}
	}
}

// A participant's fixed request headers naming a header the gateway sets
// itself keep none of them in the responder (WithBackendHeaders drops each),
// and keep a routing header configured beside them. The PA rows
// (workstream_pa_backendrequestheaders_test.go) prove no request carries one.
func TestWithBackendHeaders_KeepsNoneTheGatewaySets(t *testing.T) {
	const operators = "configured-by-the-operator"
	configured := http.Header{"X-Route-Key": {"plan-7"}}
	for _, name := range BackendRequestHeaders() {
		configured[name] = []string{operators}
	}
	n := NewNativeResponder(http.DefaultClient, "https://payer.example", nil, WithBackendHeaders(configured))
	for _, name := range BackendRequestHeaders() {
		if _, kept := n.backendHeaders[name]; kept {
			t.Errorf("WithBackendHeaders kept %s", name)
		}
	}
	if n.backendHeaders.Get("X-Route-Key") != "plan-7" {
		t.Errorf("WithBackendHeaders dropped the routing header: %v", n.backendHeaders)
	}
	// A set naming only headers the gateway sets leaves nothing to add.
	only := NewNativeResponder(http.DefaultClient, "https://payer.example", nil, WithBackendHeaders(http.Header{RequesterHeader: {operators}}))
	if only.backendHeaders != nil {
		t.Errorf("WithBackendHeaders kept %v from a set of the gateway's own headers alone", only.backendHeaders)
	}
}
