package engine

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	vocab "github.com/SmartHealthNetwork/shn-gateway/recording"
)

func TestResourceRef(t *testing.T) {
	cases := []struct {
		name    string
		in      string
		wantRef string
		wantOK  bool
	}{
		{"diagnostic report", `{"resourceType":"DiagnosticReport","id":"op-xyz","status":"final"}`, "DiagnosticReport/op-xyz", true},
		{"document reference", `{"resourceType":"DocumentReference","id":"doc-9"}`, "DocumentReference/doc-9", true},
		{"missing id", `{"resourceType":"DiagnosticReport","status":"final"}`, "", false},
		{"missing type", `{"id":"x"}`, "", false},
		{"not json", `not json`, "", false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			ref, ok := resourceRef([]byte(c.in))
			if ref != c.wantRef || ok != c.wantOK {
				t.Errorf("resourceRef = (%q,%v), want (%q,%v)", ref, ok, c.wantRef, c.wantOK)
			}
		})
	}
}

// An open order with no identity, found after the legs answered, is this
// gateway's own failure to use what its system holds: recorded other and
// marked a fault, never a refusal naming no rule. A refusal already settled
// for the call stays the call's.
func TestOrderRefOrFail_AnOrderWithNoIdentityIsTheGatewaysOwnFailure(t *testing.T) {
	for _, row := range []struct {
		name          string
		settle        func(*exchangeRecorder)
		outcome, mark string
	}{
		{"the legs answered", func(x *exchangeRecorder) { x.decided(ExchangeAnswered, "", "") }, ExchangeOther, RefusalMarkFault},
		{"a fidelity refusal settled", func(x *exchangeRecorder) { x.refusedFidelity(vocab.RefusalStageVerify) }, ExchangeRefused, RefusalFidelity},
	} {
		t.Run(row.name, func(t *testing.T) {
			x := &exchangeRecorder{self: RefusedByProviderGateway}
			x.rec.Route = "order-row"
			row.settle(x)
			rec := httptest.NewRecorder()
			ctx := context.WithValue(context.Background(), exchangeRecorderKey{}, x)
			if _, ok := orderRefOrFail(ctx, &exchangeWriter{ResponseWriter: rec, x: x}, []byte(`{"resourceType":"ServiceRequest"}`)); ok {
				t.Fatal("an order with no identity was named")
			}
			s, _, _ := x.settledFor(http.StatusBadGateway)
			if rec.Code != http.StatusBadGateway || s.outcome != row.outcome {
				t.Fatalf("answer %d settled %+v, want 502 %s", rec.Code, s, row.outcome)
			}
			if m := rec.Header().Values(RefusalHeader); len(m) != 1 || m[0] != row.mark {
				t.Fatalf("marked %q, want %q", m, row.mark)
			}
		})
	}
}
