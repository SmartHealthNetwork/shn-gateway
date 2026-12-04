package fhirsor_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"slices"
	"sync"
	"testing"

	"github.com/SmartHealthNetwork/shn-gateway/connectors/fhirsor"
	"github.com/SmartHealthNetwork/shn-gateway/internal/fhirclient"
)

// A read of the participant's system of record made under the leg's
// statement of its sender (fhirclient.WithRequester) carries it, in exactly
// one fhirclient.RequesterHeader, at the system's own origin; a redirect to
// another origin is followed with no header but Accept, Accept-Language and
// User-Agent, so the statement reaches no other origin; and a read made under
// none carries none.
func TestSoR_ARequesterStatementReachesTheSystemAlone(t *testing.T) {
	const stated = `provider-x; identifiers="http://hl7.org/fhir/sid/us-npi|1234567893"`
	var mu sync.Mutex
	var system, other []http.Header
	away := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		other = append(other, r.Header.Clone())
		mu.Unlock()
		w.Header().Set("Content-Type", "application/fhir+json")
		_, _ = w.Write([]byte(`{"resourceType":"Organization","id":"o-2"}`))
	}))
	t.Cleanup(away.Close)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		system = append(system, r.Header.Clone())
		mu.Unlock()
		if r.URL.Path == "/Organization/o-2" {
			http.Redirect(w, r, away.URL+"/Organization/o-2", http.StatusFound)
			return
		}
		w.Header().Set("Content-Type", "application/fhir+json")
		_, _ = w.Write([]byte(`{"resourceType":"Organization","id":"o-1"}`))
	}))
	t.Cleanup(srv.Close)
	sor := fhirsor.NewFromURL(srv.URL, srv.Client())
	ctx := fhirclient.WithRequester(context.Background(), stated)

	if _, found, err := sor.ResolveByReferenceContext(ctx, "Organization/o-1"); err != nil || !found {
		t.Fatalf("read: found %v, err %v", found, err)
	}
	if _, _, err := sor.ResolveByReferenceContext(ctx, "Organization/o-2"); err != nil {
		t.Fatalf("redirected read: %v", err)
	}
	if _, _, err := sor.ResolveByReferenceContext(context.Background(), "Organization/o-1"); err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(system) != 3 || len(other) != 1 {
		t.Fatalf("the system got %d reads and the other origin %d, want 3 and 1", len(system), len(other))
	}
	for i, h := range system[:2] {
		if v := h.Values(fhirclient.RequesterHeader); !slices.Equal(v, []string{stated}) {
			t.Errorf("read %d at the system carried %q, want exactly %q", i, v, stated)
		}
	}
	if v := system[2].Values(fhirclient.RequesterHeader); len(v) != 0 {
		t.Errorf("a read made under no statement carried %q", v)
	}
	if v := other[0].Values(fhirclient.RequesterHeader); len(v) != 0 {
		t.Errorf("the hop to another origin carried %q", v)
	}
}
