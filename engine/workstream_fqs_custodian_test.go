//go:build !shn_coreonly

package engine

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
)

// A federated query's token that names a custodian discloses only that
// custodian's records. The Hub routes such a token only to its custodian; a
// facility's gateway holds it to the same rule, on per-leg authority
// at every level, before it asks the consent service or reads a record. A
// token naming this facility, or naming no custodian, is answered as before.
func TestFederatedQuery_TokenNamingAnotherCustodianIsRefusedAtEveryLevel(t *testing.T) {
	t.Parallel()
	for _, level := range allLevels {
		t.Run(level.String(), func(t *testing.T) {
			p, got := newRecordingLevelPayer(t, level)
			p.answering(t, "federated-query")
			consent := &consentCounter{}
			p.g.cfg.ConsentURL = "http://consent.test"
			p.g.cfg.Client = &http.Client{Transport: consent.permits(p.g.cfg.Client.Transport)}
			reads := &lookupCounter{recordReadCounter: &recordReadCounter{SystemOfRecord: p.g.cfg.SoR, ContextSystemOfRecord: ReadSystemOfRecord(p.g.cfg.SoR)}}
			p.g.cfg.SoR = reads

			// The controls: a token naming this facility, and one naming no
			// custodian, pass to the consent check and the records, and are
			// answered from them: this payer holds none of the named type, so
			// its answer is 404 named records not held, the answer a query
			// gets once every check has passed.
			for _, custodian := range []string{p.g.cfg.HolderID, ""} {
				consent.n.Store(0)
				reads.n.Store(0)
				reads.lookups.Store(0)
				got.reset()
				ans := sendConsentedFor(t, p, "federated-query", cdexTaskFor(t, dtrFrameMember), p.pci, "Consent/c-1", custodian)
				if ans.status != http.StatusNotFound || !bytes.Contains(ans.body, []byte("named records not held")) ||
					reads.lookups.Load() == 0 || consent.n.Load() != 1 || reads.n.Load() == 0 {
					t.Fatalf("custodian %q: answer %d %s after %d patient lookups, %d consent checks and %d record reads, want 404 named records not held after the patient looked up, the consent checked once and the records read",
						custodian, ans.status, ans.body, reads.lookups.Load(), consent.n.Load(), reads.n.Load())
				}
			}

			consent.n.Store(0)
			reads.n.Store(0)
			reads.lookups.Store(0)
			got.reset()
			ans := sendConsentedFor(t, p, "federated-query", cdexTaskFor(t, dtrFrameMember), p.pci, "Consent/c-1", "another-facility")
			p.wantRefused(t, ans, http.StatusForbidden, refusalCustodianNotRecipient)
			wantRefusal(t, got.only(t), http.StatusForbidden, partyAnswering("federated-query"), RefusalAuthority)
			if n := consent.n.Load(); n != 0 {
				t.Fatalf("the facility asked the consent service %d times for a token naming another custodian", n)
			}
			if n := reads.lookups.Load(); n != 0 {
				t.Fatalf("the facility looked the patient up %d times for a token naming another custodian", n)
			}
			if n := reads.n.Load(); n != 0 {
				t.Fatalf("the facility read records %d times for a token naming another custodian", n)
			}
		})
	}
}

// lookupCounter is recordReadCounter that also counts the patient lookups,
// the first read of the system of record a federated query makes.
type lookupCounter struct {
	*recordReadCounter
	lookups atomic.Int32
}

func (c *lookupCounter) ResolvePatientContext(ctx context.Context, key string) (string, Demo, bool, error) {
	c.lookups.Add(1)
	return c.recordReadCounter.ResolvePatientContext(ctx, key)
}

// consentCounter is consentPermits that counts the consent checks it answers.
type consentCounter struct{ n atomic.Int32 }

func (c *consentCounter) permits(inner http.RoundTripper) http.RoundTripper {
	return roundTripFunc(func(r *http.Request) (*http.Response, error) {
		if r.URL.Host != "consent.test" {
			return inner.RoundTrip(r)
		}
		c.n.Add(1)
		return &http.Response{StatusCode: http.StatusOK, Header: http.Header{"Content-Type": {"application/json"}}, Request: r,
			Body: io.NopCloser(strings.NewReader(`{"permit":true,"consentRef":"Consent/c-1"}`))}, nil
	})
}
